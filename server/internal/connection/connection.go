// Package connection implements shared connection metadata and write-only secrets.
//
// Secrets are write-only and never echoed back: the API exposes only
// secret_configured / secret_version. Plaintext is used solely for server-side
// injection (execution, deployment) and never appears in responses, events,
// errors or logs.
package connection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/vault"
)

// RequestMeta carries request identifiers for auditing (shared with the identity module).
type RequestMeta = identity.RequestMeta

// Connection is externally visible connection metadata; it holds no secret values.
type Connection struct {
	ID               string         `json:"id"`
	Kind             string         `json:"kind"`
	Name             string         `json:"name"`
	Endpoint         string         `json:"endpoint"`
	Config           map[string]any `json:"config"`
	SecretConfigured bool           `json:"secret_configured"`
	SecretVersion    int            `json:"secret_version"`
	Version          int            `json:"version"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// Write is the input for creating a connection.
type Write struct {
	Kind     string         `json:"kind"`
	Name     string         `json:"name"`
	Endpoint string         `json:"endpoint"`
	Config   map[string]any `json:"config"`
	Secret   string         `json:"secret"`
}

// Update is the input for modifying a connection; SecretOperation is keep/set/clear.
type Update struct {
	Name            *string        `json:"name"`
	Endpoint        *string        `json:"endpoint"`
	Config          map[string]any `json:"config"`
	SecretOperation string         `json:"secret_operation"`
	Secret          string         `json:"secret"`
}

// Service is the single entry point for connections and secret versions.
type Service struct {
	pool  *pgxpool.Pool
	vault *vault.Vault
	now   func() time.Time
}

// New constructs the connection service. A nil vault rejects secret writes so plaintext is never silently stored without a configured key.
func New(pool *pgxpool.Pool, store *vault.Vault) *Service {
	return &Service{pool: pool, vault: store, now: func() time.Time { return time.Now().UTC() }}
}

var allowedKinds = map[string]bool{"git": true, "registry": true, "mcp": true, "smtp": true}

// List returns the active connections (metadata) in a workspace.
func (s *Service) List(ctx context.Context, workspaceID string) ([]Connection, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.kind, c.name, c.endpoint, c.config, c.version, c.created_at, c.updated_at,
		       s.id IS NOT NULL AS secret_configured,
		       coalesce(s.secret_version, 0) AS secret_version
		FROM connections c LEFT JOIN secrets s ON s.id = c.secret_id AND s.cleared_at IS NULL
		WHERE c.workspace_id = $1 AND c.deleted_at IS NULL
		ORDER BY c.created_at`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Connection, 0)
	for rows.Next() {
		item, err := scanConnection(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// Create creates a connection; secret is write-only.
func (s *Service) Create(ctx context.Context, workspaceID, actorID string, in Write, meta RequestMeta) (Connection, error) {
	if err := validateWrite(in); err != nil {
		return Connection{}, err
	}
	if in.Secret != "" && s.vault == nil {
		return Connection{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Connection{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var secretID any
	if in.Secret != "" {
		id, err := s.storeSecret(ctx, tx, workspaceID, in.Kind, in.Name, in.Secret, 1)
		if err != nil {
			return Connection{}, err
		}
		secretID = id
	}
	configJSON, err := json.Marshal(normalizeConfig(in.Config))
	if err != nil {
		return Connection{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config"})
	}
	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO connections (workspace_id, kind, name, endpoint, config, secret_id, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
		workspaceID, in.Kind, strings.TrimSpace(in.Name), strings.TrimSpace(in.Endpoint),
		configJSON, secretID, actorID).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Connection{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "connection_name_exists"})
		}
		return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.connection.create", TargetKind: "connection", TargetID: id,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"kind": in.Kind, "secret_set": in.Secret != ""},
	}); err != nil {
		return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.get(ctx, workspaceID, id)
}

// Update modifies connection metadata and the secret; masked values are never treated as a new secret.
func (s *Service) Update(ctx context.Context, workspaceID, actorID, connectionID string, in Update, ifMatch *int, meta RequestMeta) (Connection, error) {
	switch in.SecretOperation {
	case "keep", "set", "clear":
	default:
		return Connection{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "secret_operation"})
	}
	if in.SecretOperation == "set" {
		if strings.TrimSpace(in.Secret) == "" {
			return Connection{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "secret", "reason": "required"})
		}
		if IsMaskedSecret(in.Secret) {
			return Connection{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "secret", "reason": "masked_value",
			})
		}
		if s.vault == nil {
			return Connection{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Connection{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentVersion int
	var kind, name, endpoint string
	var configJSON []byte
	var currentSecretID *string
	var currentSecretVersion int
	err = tx.QueryRow(ctx, `
		SELECT c.version, c.kind, c.name, c.endpoint, c.config, c.secret_id::text,
		       coalesce(s.secret_version, 0)
		FROM connections c LEFT JOIN secrets s ON s.id = c.secret_id
		WHERE c.workspace_id = $1 AND c.id = $2 AND c.deleted_at IS NULL
		FOR UPDATE OF c`, workspaceID, connectionID,
	).Scan(&currentVersion, &kind, &name, &endpoint, &configJSON, &currentSecretID, &currentSecretVersion)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Connection{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if ifMatch != nil && *ifMatch != currentVersion {
		return Connection{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": currentVersion, "actual": *ifMatch,
		})
	}
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
		if name == "" || len([]rune(name)) > 80 {
			return Connection{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
		}
	}
	if in.Endpoint != nil {
		endpoint = strings.TrimSpace(*in.Endpoint)
		if len(endpoint) > 2048 {
			return Connection{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "endpoint"})
		}
	}
	var configValue any = configJSON
	if in.Config != nil {
		configValue, err = json.Marshal(normalizeConfig(in.Config))
		if err != nil {
			return Connection{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config"})
		}
	}

	switch in.SecretOperation {
	case "set":
		version := currentSecretVersion + 1
		id, err := s.storeSecret(ctx, tx, workspaceID, kind, name, in.Secret, version)
		if err != nil {
			return Connection{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE connections SET secret_id = $2 WHERE id = $1`, connectionID, id); err != nil {
			return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if currentSecretID != nil {
			if _, err := tx.Exec(ctx,
				`UPDATE secrets SET cleared_at = coalesce(cleared_at, now()), updated_at = now()
				 WHERE workspace_id = $1 AND id = $2`, workspaceID, *currentSecretID); err != nil {
				return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
	case "clear":
		if _, err := tx.Exec(ctx, `UPDATE connections SET secret_id = NULL WHERE id = $1`, connectionID); err != nil {
			return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if currentSecretID != nil {
			if _, err := tx.Exec(ctx,
				`UPDATE secrets SET cleared_at = now(), updated_at = now() WHERE id = $1`, *currentSecretID); err != nil {
				return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE connections SET name = $2, endpoint = $3, config = $4,
		       version = version + 1, updated_at = now()
		WHERE id = $1`, connectionID, name, endpoint, configValue); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Connection{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "connection_name_exists"})
		}
		return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.connection.update", TargetKind: "connection", TargetID: connectionID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"secret_operation": in.SecretOperation},
	}); err != nil {
		return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.get(ctx, workspaceID, connectionID)
}

// Delete removes a connection and clears its secret versions after verifying no active resources reference it.
func (s *Service) Delete(ctx context.Context, workspaceID, actorID, connectionID string, meta RequestMeta) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var secretID *string
	err = tx.QueryRow(ctx, `
		SELECT secret_id::text FROM connections
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, connectionID).Scan(&secretID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := s.checkConnectionReferencesTx(ctx, tx, workspaceID, connectionID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE connections SET deleted_at = now(), version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, connectionID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if secretID != nil {
		if _, err := tx.Exec(ctx,
			`UPDATE secrets SET cleared_at = coalesce(cleared_at, now()), updated_at = now()
			 WHERE workspace_id = $1 AND id = $2`, workspaceID, *secretID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.connection.delete", TargetKind: "connection", TargetID: connectionID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// checkConnectionReferencesTx rejects deletion while any active app, latest app environment config, or agent references the connection.
func (s *Service) checkConnectionReferencesTx(ctx context.Context, tx pgx.Tx, workspaceID, connectionID string) error {
	var appCount, configCount, agentCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM apps
		WHERE workspace_id = $1 AND deleted_at IS NULL
		  AND (
			source_connection_id = $2
			OR source_config->>'connection_id' = $2::text
			OR source_config->>'registry_connection_id' = $2::text
		  )`, workspaceID, connectionID).Scan(&appCount); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.QueryRow(ctx, `
		SELECT count(DISTINCT a.id)
		FROM apps a
		JOIN (
			SELECT DISTINCT ON (app_id, environment_id) app_id, environment_id, topology
			FROM app_env_configs
			WHERE workspace_id = $1
			ORDER BY app_id, environment_id, config_version DESC
		) latest ON latest.app_id = a.id
		CROSS JOIN LATERAL jsonb_array_elements(
			CASE WHEN jsonb_typeof(latest.topology->'components') = 'array'
			     THEN latest.topology->'components' ELSE '[]'::jsonb END
		) comp
		WHERE a.workspace_id = $1 AND a.deleted_at IS NULL
		  AND comp->>'registry_connection_id' = $2::text`,
		workspaceID, connectionID).Scan(&configCount); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.QueryRow(ctx, `
		SELECT count(DISTINCT a.id)
		FROM agents a
		JOIN agent_config_versions c
		  ON c.workspace_id = a.workspace_id AND c.agent_id = a.id AND c.version = a.config_version
		CROSS JOIN LATERAL jsonb_array_elements(
			CASE WHEN jsonb_typeof(c.mcp_servers) = 'array'
			     THEN c.mcp_servers ELSE '[]'::jsonb END
		) mcp
		WHERE a.workspace_id = $1 AND a.deleted_at IS NULL
		  AND mcp->>'connection_id' = $2::text`,
		workspaceID, connectionID).Scan(&agentCount); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if appCount > 0 || configCount > 0 || agentCount > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason":           "connection_in_use",
			"apps":             appCount,
			"app_env_configs":  configCount,
			"agents":           agentCount,
		})
	}
	return nil
}

// ResolveSecret is only called for server-internal injection; it returns plaintext, which callers must never log or return in a response.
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
		if errors.Is(err, pgx.ErrNoRows) {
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

func (s *Service) get(ctx context.Context, workspaceID, connectionID string) (Connection, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT c.id, c.kind, c.name, c.endpoint, c.config, c.version, c.created_at, c.updated_at,
		       s.id IS NOT NULL AS secret_configured,
		       coalesce(s.secret_version, 0) AS secret_version
		FROM connections c LEFT JOIN secrets s ON s.id = c.secret_id AND s.cleared_at IS NULL
		WHERE c.workspace_id = $1 AND c.id = $2 AND c.deleted_at IS NULL`, workspaceID, connectionID)
	item, err := scanConnection(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Connection{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Connection{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return item, nil
}

type scanner interface{ Scan(dest ...any) error }

func scanConnection(row scanner) (Connection, error) {
	var item Connection
	var configJSON []byte
	if err := row.Scan(&item.ID, &item.Kind, &item.Name, &item.Endpoint, &configJSON,
		&item.Version, &item.CreatedAt, &item.UpdatedAt, &item.SecretConfigured, &item.SecretVersion); err != nil {
		return Connection{}, err
	}
	item.Config = decodeConfig(configJSON)
	return item, nil
}

func (s *Service) storeSecret(ctx context.Context, tx pgx.Tx, workspaceID, kind, name, secret string, version int) (string, error) {
	if IsMaskedSecret(secret) {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "secret", "reason": "masked_value"})
	}
	sealed, err := s.vault.Seal([]byte(secret))
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	// key_hint is for human identification only and contains no key material.
	hint := kind + ":" + name
	if len(hint) > 120 {
		hint = hint[:120]
	}
	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1, 'connection', $2, $3, $4, $5) RETURNING id`,
		workspaceID, hint, sealed, s.vault.Version(), version).Scan(&id)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	return id, nil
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
	out := map[string]any{}
	if len(raw) == 0 {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}
