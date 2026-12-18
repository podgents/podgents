package app

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type connectionRow struct {
	endpoint string
	config   []byte
	secretID *string
}

func parseConnectionEndpoint(r connectionRow) (host, username string) {
	host = r.endpoint
	if len(r.config) > 0 {
		settings := map[string]any{}
		if json.Unmarshal(r.config, &settings) == nil {
			if value, ok := settings["username"].(string); ok {
				username = value
			}
			if value, ok := settings["host"].(string); ok && value != "" {
				host = value
			}
		}
	}
	return host, username
}

func (s *Service) loadConnectionAuth(ctx context.Context, q sqlkit.Querier, workspaceID, connectionID, kind, field string) (*BuildAuth, string, error) {
	if connectionID == "" {
		return nil, "", nil
	}
	var r connectionRow
	err := q.QueryRow(ctx, `
		SELECT endpoint, config, secret_id::text FROM connections
		WHERE workspace_id = $1 AND id = $2 AND kind = $3 AND deleted_at IS NULL`,
		workspaceID, connectionID, kind).Scan(&r.endpoint, &r.config, &r.secretID)
	if sqlkit.IsNotFound(err) {
		return nil, "", fmt.Errorf("%s connection is not available", field)
	}
	if err != nil {
		return nil, "", err
	}
	host, username := parseConnectionEndpoint(r)
	if host == "" {
		return nil, "", fmt.Errorf("%s connection has no endpoint", field)
	}
	if r.secretID == nil {
		return &BuildAuth{Host: host, Username: username}, host, nil
	}
	if s.vault == nil {
		return nil, "", fmt.Errorf("secret key not configured")
	}
	var ciphertext []byte
	var cleared *time.Time
	if err := q.QueryRow(ctx, `
		SELECT ciphertext, cleared_at FROM secrets
		WHERE workspace_id = $1 AND id = $2`, workspaceID, *r.secretID).Scan(&ciphertext, &cleared); err != nil {
		return nil, "", fmt.Errorf("%s connection secret is not available", field)
	}
	if cleared != nil {
		return nil, "", fmt.Errorf("%s connection secret was cleared", field)
	}
	plaintext, err := s.vault.Open(ciphertext)
	if err != nil {
		return nil, "", fmt.Errorf("%s connection secret cannot be decrypted", field)
	}
	if username == "" {
		username = defaultTokenUsername(host)
	}
	return &BuildAuth{Host: host, Username: username, Password: string(plaintext)}, host, nil
}

// RegistryPullAuths resolves registry connection credentials in memory using batched connection and secret lookups.
func (s *Service) RegistryPullAuths(ctx context.Context, workspaceID string, connectionIDs []string) (map[string]RegistryPullAuth, error) {
	ids := sqlkit.UniqueNonEmpty(connectionIDs)
	out := make(map[string]RegistryPullAuth, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	canonByRaw := make(map[string]string, len(ids))
	canonIDs := make([]string, 0, len(ids))
	for _, connectionID := range ids {
		parsed, err := uuid.Parse(connectionID)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "registry_connection_id", "reason": "invalid_uuid"})
		}
		canon := parsed.String()
		canonByRaw[connectionID] = canon
		canonIDs = append(canonIDs, canon)
	}
	canonIDs = sqlkit.UniqueNonEmpty(canonIDs)
	conns, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT id::text, endpoint, config, secret_id::text FROM connections
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND kind = 'registry' AND deleted_at IS NULL`,
		func(row sqlkit.Scanner) (string, connectionRow, error) {
			var id string
			var r connectionRow
			err := row.Scan(&id, &r.endpoint, &r.config, &r.secretID)
			return id, r, err
		}, workspaceID, canonIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "registry_credential_unavailable", "connection_id": ids[0], "detail": err.Error(),
		})
	}
	secretIDs := make([]string, 0, len(conns))
	for _, r := range conns {
		if r.secretID != nil && *r.secretID != "" {
			secretIDs = append(secretIDs, *r.secretID)
		}
	}
	type secretCipher struct {
		ciphertext []byte
		cleared    *time.Time
	}
	secrets := map[string]secretCipher{}
	var secretLoadErr error
	if uniqueSecretIDs := sqlkit.UniqueNonEmpty(secretIDs); len(uniqueSecretIDs) > 0 && s.vault != nil {
		loaded, sErr := sqlkit.QueryMap(ctx, s.pool, `
			SELECT id::text, ciphertext, cleared_at FROM secrets
			WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
			func(row sqlkit.Scanner) (string, secretCipher, error) {
				var id string
				var sc secretCipher
				err := row.Scan(&id, &sc.ciphertext, &sc.cleared)
				return id, sc, err
			}, workspaceID, uniqueSecretIDs)
		if sErr != nil {
			secretLoadErr = sErr
		} else {
			secrets = loaded
		}
	}
	credErr := func(connectionID, detail string) error {
		return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "registry_credential_unavailable", "connection_id": connectionID, "detail": detail,
		})
	}
	for _, connectionID := range ids {
		r, ok := conns[canonByRaw[connectionID]]
		if !ok {
			return nil, credErr(connectionID, "registry connection is not available")
		}
		host, username := parseConnectionEndpoint(r)
		if host == "" {
			return nil, credErr(connectionID, "registry connection has no endpoint")
		}
		if r.secretID == nil {
			out[connectionID] = RegistryPullAuth{ConnectionID: connectionID, Host: host, Username: username}
			continue
		}
		if s.vault == nil {
			return nil, credErr(connectionID, "secret key not configured")
		}
		if secretLoadErr != nil {
			return nil, credErr(connectionID, secretLoadErr.Error())
		}
		sc, ok := secrets[*r.secretID]
		if !ok {
			return nil, credErr(connectionID, "registry connection secret is not available")
		}
		if sc.cleared != nil {
			return nil, credErr(connectionID, "registry connection secret was cleared")
		}
		plaintext, err := s.vault.Open(sc.ciphertext)
		if err != nil {
			return nil, credErr(connectionID, "registry connection secret cannot be decrypted")
		}
		if username == "" {
			username = defaultTokenUsername(host)
		}
		out[connectionID] = RegistryPullAuth{
			ConnectionID: connectionID, Host: host, Username: username, Password: string(plaintext),
		}
	}
	return out, nil
}

func (s *Service) resolveBuildCredentials(ctx context.Context, tx pgx.Tx, workspaceID string,
	params *BuildParams) (*BuildAuth, *BuildAuth, error) {
	if params.Git != nil {
		gitAuth, _, err := s.loadConnectionAuth(ctx, tx, workspaceID, params.Git.ConnectionID, "git", "git")
		if err != nil {
			return nil, nil, err
		}
		var registryAuth *BuildAuth
		if params.Git.RegistryConnectionID != "" {
			auth, host, err := s.loadConnectionAuth(ctx, tx, workspaceID, params.Git.RegistryConnectionID, "registry", "registry")
			if err != nil {
				return nil, nil, err
			}
			if auth != nil && auth.Host == "" {
				auth.Host = host
			}
			registryAuth = auth
		}
		return gitAuth, registryAuth, nil
	}
	if params.Image != nil {
		auth, _, err := s.loadConnectionAuth(ctx, tx, workspaceID, params.Image.ConnectionID, "registry", "registry")
		if err != nil {
			return nil, nil, err
		}
		return nil, auth, nil
	}
	return nil, nil, nil
}
