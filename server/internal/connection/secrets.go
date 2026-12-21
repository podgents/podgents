package connection

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

var allowedKinds = map[string]bool{"git": true, "registry": true, "mcp": true, "smtp": true}

// ResolveSecret returns plaintext for server-internal injection; callers must never log or echo it.
func (s *Service) ResolveSecret(ctx context.Context, workspaceID, secretID string) (string, error) {
	if s.vault == nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	var ciphertext []byte
	var clearedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT ciphertext, cleared_at FROM secrets
		WHERE workspace_id = $1 AND id = $2`, workspaceID, secretID).Scan(&ciphertext, &clearedAt)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return "", v1.NewAPIError(v1.ErrSecretRefUnavailable, nil)
		}
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	if clearedAt != nil {
		return "", v1.NewAPIError(v1.ErrSecretRefUnavailable, nil)
	}
	plaintext, err := s.vault.Open(ciphertext)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrSecretRefUnavailable, nil)
	}
	return string(plaintext), nil
}

func (s *Service) storeSecret(ctx context.Context, tx pgx.Tx, workspaceID, kind, name, secret string, version int) (string, error) {
	if IsMaskedSecret(secret) {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "secret", "reason": "masked_value"})
	}
	sealed, err := s.vault.Seal([]byte(secret))
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	hint := kind + ":" + name
	if len(hint) > 120 {
		hint = hint[:120]
	}
	id, err := sqlkit.QueryScalar[string](ctx, tx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1, 'connection', $2, $3, $4, $5) RETURNING id`,
		workspaceID, hint, sealed, s.vault.Version(), version)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	return id, nil
}

func (s *Service) validateSecretOperation(in Update) error {
	switch in.SecretOperation {
	case "keep", "set", "clear":
	default:
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "secret_operation"})
	}
	if in.SecretOperation != "set" {
		return nil
	}
	if strings.TrimSpace(in.Secret) == "" {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "secret", "reason": "required"})
	}
	if IsMaskedSecret(in.Secret) {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "secret", "reason": "masked_value"})
	}
	if s.vault == nil {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	return nil
}

func validateWrite(in Write) error {
	if !allowedKinds[in.Kind] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "kind"})
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 80 {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	if len(strings.TrimSpace(in.Endpoint)) > 2048 {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "endpoint"})
	}
	if IsMaskedSecret(in.Secret) {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "secret", "reason": "masked_value"})
	}
	return nil
}

// IsMaskedSecret detects masked values echoed back by the UI so a mask is never stored as a new secret.
func IsMaskedSecret(value string) bool {
	value = strings.TrimSpace(value)
	if len([]rune(value)) < 4 {
		return false
	}
	for _, r := range value {
		switch r {
		case '•', '*', '·', '●':
		default:
			return false
		}
	}
	return true
}

func normalizeConfig(config map[string]any) map[string]any {
	if config == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(config))
	for key, value := range config {
		key = strings.TrimSpace(key)
		if key == "" || isSensitiveKey(key) {
			continue
		}
		out[key] = value
	}
	return out
}

func isSensitiveKey(key string) bool {
	lower := strings.ToLower(key)
	for _, token := range []string{"secret", "password", "token", "private_key", "credential"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func decodeConfig(raw []byte) map[string]any {
	out := sqlkit.UnmarshalJSONOr[map[string]any](raw, nil)
	if out == nil {
		return map[string]any{}
	}
	return out
}
