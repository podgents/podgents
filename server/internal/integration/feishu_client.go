package integration

import (
	"context"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) loadIntegrationWithSecrets(ctx context.Context, workspaceID, agentID, integrationID string) (integrationRow, map[string]string, error) {
	if _, err := uuid.Parse(integrationID); err != nil {
		return integrationRow{}, nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return s.loadRuntimeIntegrationAndSecrets(ctx, `
		SELECT `+integrationRuntimeColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.id = $3`, workspaceID, agentID, integrationID)
}

func (s *Service) loadIntegrationByPathToken(ctx context.Context, provider, pathToken string) (integrationRow, map[string]string, error) {
	return s.loadRuntimeIntegrationAndSecrets(ctx, `
		SELECT `+integrationRuntimeColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
		WHERE i.provider = $1 AND i.path_token = $2`, provider, strings.TrimSpace(pathToken))
}

func (s *Service) loadIntegrationByID(ctx context.Context, integrationID string) (integrationRow, map[string]string, error) {
	return s.loadRuntimeIntegrationAndSecrets(ctx, `
		SELECT `+integrationRuntimeColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
		WHERE i.id = $1`, integrationID)
}

func (s *Service) loadRuntimeIntegrationAndSecrets(ctx context.Context, query string, args ...any) (integrationRow, map[string]string, error) {
	row, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), query, scanIntegrationRow, args...)
	if err != nil {
		return integrationRow{}, nil, mapQueryError(err)
	}
	secrets, err := s.openSecretMap(ctx, s.pool, row.WorkspaceID, row.SecretID, "agent_integration")
	if err != nil {
		return integrationRow{}, nil, err
	}
	return row, secrets, nil
}

// loadIntegrationsWithSecretsByIDs batch-loads active integrations and their secrets in two queries.
func (s *Service) loadIntegrationsWithSecretsByIDs(ctx context.Context, integrationIDs []string) map[string]loadedIntegration {
	ids := sqlkit.UniqueNonEmpty(integrationIDs)
	if len(ids) == 0 {
		return nil
	}
	rows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+integrationRuntimeColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
		WHERE i.id = ANY($1::uuid[]) AND i.enabled = true`, scanIntegrationRow, ids)
	if err != nil || len(rows) == 0 {
		return nil
	}
	secretIDs := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.SecretID != "" {
			secretIDs = append(secretIDs, r.SecretID)
		}
	}
	sealed := s.loadSealedSecretsByIDs(ctx, secretIDs, "agent_integration")
	out := make(map[string]loadedIntegration, len(rows))
	for _, r := range rows {
		secrets, err := s.unsealRowSecret(r.WorkspaceID, r.SecretID, sealed)
		if err != nil {
			continue
		}
		out[r.ID] = loadedIntegration{row: r, secrets: secrets}
	}
	return out
}

func (s *Service) newFeishuClient(appID, appSecret, region string) *feishu.Client {
	return feishu.NewClient(appID, appSecret, feishu.ClientOptions{
		Region:     feishu.NormalizeRegion(region),
		BaseURL:    s.feishuBaseURL,
		HTTPClient: s.httpClient,
	})
}

func (s *Service) clientForRow(row integrationRow, secrets map[string]string) *feishu.Client {
	appID := stringVal(row.Config, "app_id")
	region := feishu.NormalizeRegion(stringVal(row.Config, "region"))
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if cached, ok := s.clients[row.ID]; ok && cached.appID == appID && cached.region == region && cached.secretVersion == row.SecretVersion {
		return cached.client
	}
	client := s.newFeishuClient(appID, secrets["app_secret"], region)
	s.clients[row.ID] = &cachedFeishuClient{
		appID:         appID,
		region:        region,
		secretVersion: row.SecretVersion,
		client:        client,
	}
	return client
}

func (s *Service) dropCachedClient(integrationID string) {
	s.clientMu.Lock()
	delete(s.clients, integrationID)
	s.clientMu.Unlock()
}
