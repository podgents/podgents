package infra

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// DNSCredential is metadata for a workspace DNS-01 provider credential.
// Secret values are write-only and never echoed in responses.
type DNSCredential struct {
	ID                    string    `json:"id"`
	Name                  string    `json:"name"`
	Provider              string    `json:"provider"`
	Configured            bool      `json:"configured"`
	BoundCertificateCount int       `json:"bound_certificate_count"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

// DNSCredentialInput is the request to create a workspace DNS credential.
type DNSCredentialInput struct {
	Name        string            `json:"name"`
	Provider    string            `json:"provider"`
	Credentials map[string]string `json:"credentials"`
}

// DNSCredentialUpdateInput is the request to rename or rotate a DNS credential.
type DNSCredentialUpdateInput struct {
	Name        *string           `json:"name,omitempty"`
	Credentials map[string]string `json:"credentials,omitempty"`
}

// ListDNSCredentials returns metadata for all active DNS provider credentials in a workspace.
func (s *Service) ListDNSCredentials(ctx context.Context, workspaceID string) ([]DNSCredential, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT d.id::text, d.name, d.provider, (s.id IS NOT NULL) AS configured,
		       coalesce((SELECT count(*) FROM certificates c WHERE c.dns_credential_id = d.id AND c.deleted_at IS NULL), 0),
		       d.created_at, d.updated_at
		FROM dns_credentials d
		LEFT JOIN secrets s ON s.id = d.secret_id AND s.cleared_at IS NULL
		WHERE d.workspace_id = $1 AND d.deleted_at IS NULL
		ORDER BY d.created_at DESC`, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]DNSCredential, 0)
	for rows.Next() {
		var item DNSCredential
		if err := rows.Scan(&item.ID, &item.Name, &item.Provider, &item.Configured,
			&item.BoundCertificateCount, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, errUnavailable("")
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// GetDNSCredential returns metadata for one workspace DNS credential.
func (s *Service) GetDNSCredential(ctx context.Context, workspaceID, credentialID string) (DNSCredential, error) {
	if !isUUID(credentialID) {
		return DNSCredential{}, errInvalid("credential_id", "")
	}
	var item DNSCredential
	err := s.pool.QueryRow(ctx, `
		SELECT d.id::text, d.name, d.provider, (s.id IS NOT NULL) AS configured,
		       coalesce((SELECT count(*) FROM certificates c WHERE c.dns_credential_id = d.id AND c.deleted_at IS NULL), 0),
		       d.created_at, d.updated_at
		FROM dns_credentials d
		LEFT JOIN secrets s ON s.id = d.secret_id AND s.cleared_at IS NULL
		WHERE d.workspace_id = $1 AND d.id = $2 AND d.deleted_at IS NULL`,
		workspaceID, credentialID).Scan(&item.ID, &item.Name, &item.Provider, &item.Configured,
		&item.BoundCertificateCount, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DNSCredential{}, errNotFound()
		}
		return DNSCredential{}, errUnavailable("")
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

// CreateDNSCredential validates, encrypts, and stores a workspace DNS provider credential.
func (s *Service) CreateDNSCredential(ctx context.Context, workspaceID, actorID string, in DNSCredentialInput, meta RequestMeta) (DNSCredential, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return DNSCredential{}, errInvalid("name", "required")
	}
	if len([]rune(name)) > 120 {
		return DNSCredential{}, errInvalid("name", "too_long")
	}
	provider, cleaned, err := validateDNSProviderCredentials(in.Provider, in.Credentials)
	if err != nil {
		return DNSCredential{}, err
	}
	if s.vault == nil {
		return DNSCredential{}, errSecretUnavailable()
	}
	secretPayload, err := json.Marshal(cleaned)
	if err != nil {
		return DNSCredential{}, errUnavailable("")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return DNSCredential{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra.dns_credential", provider, string(secretPayload))
	if err != nil {
		return DNSCredential{}, err
	}
	now := s.now()
	var credentialID string
	err = tx.QueryRow(ctx, `
		INSERT INTO dns_credentials (workspace_id, name, provider, secret_id, created_by, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`,
		workspaceID, name, provider, secretID, actorID, now).Scan(&credentialID)
	if err != nil {
		if sqlkit.IsUniqueViolation(err) {
			return DNSCredential{}, errConflict("dns_credential_name_taken", map[string]any{"name": name})
		}
		return DNSCredential{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.dns_credential.create", TargetKind: "dns_credential", TargetID: credentialID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"name": name, "provider": provider, "detail": "凭据只写，未记录明文",
		},
	}); err != nil {
		return DNSCredential{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return DNSCredential{}, errUnavailable("")
	}
	return s.GetDNSCredential(ctx, workspaceID, credentialID)
}

// UpdateDNSCredential updates the name and/or rotates the encrypted secret of a DNS credential.
func (s *Service) UpdateDNSCredential(ctx context.Context, workspaceID, credentialID, actorID string, in DNSCredentialUpdateInput, meta RequestMeta) (DNSCredential, error) {
	if !isUUID(credentialID) {
		return DNSCredential{}, errInvalid("credential_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return DNSCredential{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentName, provider, oldSecretID string
	if err := tx.QueryRow(ctx, `
		SELECT name, provider, secret_id::text
		FROM dns_credentials
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
		workspaceID, credentialID).Scan(&currentName, &provider, &oldSecretID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DNSCredential{}, errNotFound()
		}
		return DNSCredential{}, errUnavailable("")
	}

	nextName := currentName
	if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
		if trimmed == "" {
			return DNSCredential{}, errInvalid("name", "required")
		}
		if len([]rune(trimmed)) > 120 {
			return DNSCredential{}, errInvalid("name", "too_long")
		}
		nextName = trimmed
	}

	nextSecretID := oldSecretID
	rotated := false
	if len(in.Credentials) > 0 {
		if s.vault == nil {
			return DNSCredential{}, errSecretUnavailable()
		}
		_, cleaned, err := validateDNSProviderCredentials(provider, in.Credentials)
		if err != nil {
			return DNSCredential{}, err
		}
		payload, err := json.Marshal(cleaned)
		if err != nil {
			return DNSCredential{}, errUnavailable("")
		}
		nextSecretID, err = s.storeSecretTx(ctx, tx, workspaceID, "infra.dns_credential", provider, string(payload))
		if err != nil {
			return DNSCredential{}, err
		}
		rotated = true
	}

	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE dns_credentials SET name = $3, secret_id = $4, updated_at = $5
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, credentialID, nextName, nextSecretID, now); err != nil {
		if sqlkit.IsUniqueViolation(err) {
			return DNSCredential{}, errConflict("dns_credential_name_taken", map[string]any{"name": nextName})
		}
		return DNSCredential{}, errUnavailable("")
	}
	if rotated && oldSecretID != "" && oldSecretID != nextSecretID {
		if _, err := tx.Exec(ctx, `
			UPDATE secrets SET cleared_at = $2 WHERE workspace_id = $1 AND id = $3 AND cleared_at IS NULL`,
			workspaceID, now, oldSecretID); err != nil {
			return DNSCredential{}, errUnavailable("")
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.dns_credential.update", TargetKind: "dns_credential", TargetID: credentialID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": nextName, "provider": provider, "rotated": rotated},
	}); err != nil {
		return DNSCredential{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return DNSCredential{}, errUnavailable("")
	}
	return s.GetDNSCredential(ctx, workspaceID, credentialID)
}

// DeleteDNSCredential soft-deletes a DNS credential and clears its encrypted secret if unused.
func (s *Service) DeleteDNSCredential(ctx context.Context, workspaceID, credentialID, actorID string, meta RequestMeta) error {
	if !isUUID(credentialID) {
		return errInvalid("credential_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var bound int
	var secretID string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce((SELECT count(*) FROM certificates c WHERE c.dns_credential_id = d.id AND c.deleted_at IS NULL), 0),
		       d.secret_id::text
		FROM dns_credentials d
		WHERE d.workspace_id = $1 AND d.id = $2 AND d.deleted_at IS NULL FOR UPDATE`,
		workspaceID, credentialID).Scan(&bound, &secretID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound()
		}
		return errUnavailable("")
	}
	if bound > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "dns_credential_in_use", "bound_certificates": bound,
			"detail": "先解除证书对 DNS 凭据的绑定或更换凭据",
		})
	}
	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE dns_credentials SET deleted_at = $2, updated_at = $2 WHERE workspace_id = $1 AND id = $3`,
		workspaceID, now, credentialID); err != nil {
		return errUnavailable("")
	}
	if secretID != "" {
		if _, err := tx.Exec(ctx, `
			UPDATE secrets SET cleared_at = $2 WHERE workspace_id = $1 AND id = $3 AND cleared_at IS NULL`,
			workspaceID, now, secretID); err != nil {
			return errUnavailable("")
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.dns_credential.delete", TargetKind: "dns_credential", TargetID: credentialID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return errUnavailable("")
	}
	return tx.Commit(ctx)
}

// buildDNSProvider decrypts a workspace DNS credential in memory and builds the matching DNSProvider.
func (s *Service) buildDNSProvider(ctx context.Context, workspaceID, credentialID string) (DNSProvider, error) {
	var provider, secretID string
	if err := s.pool.QueryRow(ctx, `
		SELECT provider, secret_id::text
		FROM dns_credentials
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, credentialID).Scan(&provider, &secretID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "dns_credential_unavailable",
				"detail": "关联的 DNS 凭据不存在或已删除",
			})
		}
		return nil, errUnavailable("")
	}
	raw, err := s.openSecret(ctx, workspaceID, secretID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "dns_credential_unavailable",
			"detail": "DNS 凭据密钥不可用",
		})
	}
	creds := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &creds); err != nil {
		return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "dns_credential_invalid",
			"detail": "DNS 凭据格式无效",
		})
	}
	factory := s.opts.DNSProviderFactory
	if factory == nil {
		factory = defaultDNSProviderFactory
	}
	return factory(provider, creds, &http.Client{Timeout: 20 * time.Second})
}
