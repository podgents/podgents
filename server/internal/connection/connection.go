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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/vault"
)

// RequestMeta carries request identifiers for auditing.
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
}

// New constructs the connection service. A nil vault rejects secret writes so plaintext is never stored.
func New(pool *pgxpool.Pool, store *vault.Vault) *Service {
	return &Service{pool: pool, vault: store}
}

const connectionSelectFrom = `
	SELECT c.id, c.kind, c.name, c.endpoint, c.config, c.version, c.created_at, c.updated_at,
	       s.id IS NOT NULL AS secret_configured,
	       coalesce(s.secret_version, 0) AS secret_version
	FROM connections c LEFT JOIN secrets s ON s.id = c.secret_id AND s.cleared_at IS NULL`

// List returns the active connections (metadata) in a workspace.
func (s *Service) List(ctx context.Context, workspaceID string) ([]Connection, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, connectionSelectFrom+`
		WHERE c.workspace_id = $1 AND c.deleted_at IS NULL
		ORDER BY c.created_at`, scanConnection, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

// Create creates a connection; secret is write-only.
func (s *Service) Create(ctx context.Context, workspaceID, actorID string, in Write, meta RequestMeta) (Connection, error) {
	if err := validateWrite(in); err != nil {
		return Connection{}, err
	}
	if in.Secret != "" && s.vault == nil {
		return Connection{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	configJSON, err := json.Marshal(normalizeConfig(in.Config))
	if err != nil {
		return Connection{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config"})
	}

	id, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		var secretID any
		if in.Secret != "" {
			sid, err := s.storeSecret(ctx, tx, workspaceID, in.Kind, in.Name, in.Secret, 1)
			if err != nil {
				return "", err
			}
			secretID = sid
		}
		connID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO connections (workspace_id, kind, name, endpoint, config, secret_id, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
			workspaceID, in.Kind, strings.TrimSpace(in.Name), strings.TrimSpace(in.Endpoint),
			configJSON, secretID, actorID)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "connection_name_exists"})
			}
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.connection.create", TargetKind: "connection", TargetID: connID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"kind": in.Kind, "secret_set": in.Secret != ""},
		}); err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		return connID, nil
	})
	if err != nil {
		return Connection{}, mapAPIError(err, v1.ErrInternal)
	}
	return s.get(ctx, workspaceID, id)
}

// Update modifies connection metadata and the secret; masked values are never treated as a new secret.
func (s *Service) Update(ctx context.Context, workspaceID, actorID, connectionID string, in Update, ifMatch *int, meta RequestMeta) (Connection, error) {
	if err := s.validateSecretOperation(in); err != nil {
		return Connection{}, err
	}

	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var currentVersion, currentSecretVersion int
		var kind, name, endpoint string
		var configJSON []byte
		var currentSecretID *string
		err := tx.QueryRow(ctx, `
			SELECT c.version, c.kind, c.name, c.endpoint, c.config, c.secret_id::text,
			       coalesce(s.secret_version, 0)
			FROM connections c LEFT JOIN secrets s ON s.id = c.secret_id
			WHERE c.workspace_id = $1 AND c.id = $2 AND c.deleted_at IS NULL
			FOR UPDATE OF c`, workspaceID, connectionID,
		).Scan(&currentVersion, &kind, &name, &endpoint, &configJSON, &currentSecretID, &currentSecretVersion)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return v1.NewAPIError(v1.ErrNotFound, nil)
			}
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if ifMatch != nil && *ifMatch != currentVersion {
			return v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": currentVersion, "actual": *ifMatch})
		}
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
			if name == "" || len([]rune(name)) > 80 {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
			}
		}
		if in.Endpoint != nil {
			endpoint = strings.TrimSpace(*in.Endpoint)
			if len(endpoint) > 2048 {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "endpoint"})
			}
		}
		var configValue any = configJSON
		if in.Config != nil {
			configValue, err = json.Marshal(normalizeConfig(in.Config))
			if err != nil {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config"})
			}
		}

		upd := sqlkit.NewUpdate("connections").
			Set("name", name).
			Set("endpoint", endpoint).
			Set("config", configValue).
			SetExpr("version = version + 1").
			SetExpr("updated_at = now()")

		switch in.SecretOperation {
		case "set":
			id, err := s.storeSecret(ctx, tx, workspaceID, kind, name, in.Secret, currentSecretVersion+1)
			if err != nil {
				return err
			}
			upd.Set("secret_id", id)
		case "clear":
			upd.SetExpr("secret_id = NULL")
		}
		upd.WhereEq("id", connectionID)

		query, args := upd.Build()
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "connection_name_exists"})
			}
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if currentSecretID != nil && (in.SecretOperation == "set" || in.SecretOperation == "clear") {
			if _, err := tx.Exec(ctx,
				`UPDATE secrets SET cleared_at = coalesce(cleared_at, now()), updated_at = now()
				 WHERE workspace_id = $1 AND id = $2`, workspaceID, *currentSecretID); err != nil {
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.connection.update", TargetKind: "connection", TargetID: connectionID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"secret_operation": in.SecretOperation},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		return Connection{}, mapAPIError(err, v1.ErrInternal)
	}
	return s.get(ctx, workspaceID, connectionID)
}

// Delete removes a connection and clears its secret versions after verifying no active resources reference it.
func (s *Service) Delete(ctx context.Context, workspaceID, actorID, connectionID string, meta RequestMeta) error {
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		secretID, err := sqlkit.QueryScalar[*string](ctx, tx, `
			SELECT secret_id::text FROM connections
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			FOR UPDATE`, workspaceID, connectionID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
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
		return nil
	})
	return mapAPIError(err, v1.ErrInternal)
}

// checkConnectionReferencesTx rejects deletion while any active app, latest app environment config, or agent references the connection.
func (s *Service) checkConnectionReferencesTx(ctx context.Context, tx pgx.Tx, workspaceID, connectionID string) error {
	var appCount, configCount, agentCount int
	if err := tx.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM apps
			 WHERE workspace_id = $1 AND deleted_at IS NULL
			   AND (
				source_connection_id = $2
				OR source_config->>'connection_id' = $2::text
				OR source_config->>'registry_connection_id' = $2::text
			   )),
			(SELECT count(DISTINCT a.id)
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
			   AND comp->>'registry_connection_id' = $2::text),
			(SELECT count(DISTINCT a.id)
			 FROM agents a
			 JOIN agent_config_versions c
			   ON c.workspace_id = a.workspace_id AND c.agent_id = a.id AND c.version = a.config_version
			 CROSS JOIN LATERAL jsonb_array_elements(
				CASE WHEN jsonb_typeof(c.mcp_servers) = 'array'
				     THEN c.mcp_servers ELSE '[]'::jsonb END
			 ) mcp
			 WHERE a.workspace_id = $1 AND a.deleted_at IS NULL
			   AND mcp->>'connection_id' = $2::text)`,
		workspaceID, connectionID).Scan(&appCount, &configCount, &agentCount); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if appCount > 0 || configCount > 0 || agentCount > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason":          "connection_in_use",
			"apps":            appCount,
			"app_env_configs": configCount,
			"agents":          agentCount,
		})
	}
	return nil
}

func (s *Service) get(ctx context.Context, workspaceID, connectionID string) (Connection, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), connectionSelectFrom+`
		WHERE c.workspace_id = $1 AND c.id = $2 AND c.deleted_at IS NULL`,
		scanConnection, workspaceID, connectionID)
	if err != nil {
		return Connection{}, mapAPIError(err, v1.ErrInternal)
	}
	return item, nil
}

func scanConnection(row sqlkit.Scanner) (Connection, error) {
	var item Connection
	var configJSON []byte
	if err := row.Scan(&item.ID, &item.Kind, &item.Name, &item.Endpoint, &configJSON,
		&item.Version, &item.CreatedAt, &item.UpdatedAt, &item.SecretConfigured, &item.SecretVersion); err != nil {
		return Connection{}, err
	}
	item.Config = decodeConfig(configJSON)
	return item, nil
}

func mapAPIError(err error, fallback v1.ErrorCode) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(v1.APIError); ok {
		return err
	}
	return v1.NewAPIError(fallback, nil)
}
