package integration

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/file"
	runsvc "github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

// Options configures optional dependencies and test overrides for Service.
type Options struct {
	Logger           *slog.Logger
	Vault            *vault.Vault
	PublicURL        string
	Now              func() time.Time
	HTTPClient       *http.Client
	FeishuBaseURL    string
	FeishuAccountURL string
}

// Service owns Agent external integrations, Feishu bidirectional messaging,
// external identity bindings, and personal push notification channels.
type Service struct {
	pool             *pgxpool.Pool
	agents           *agent.Service
	topics           *topic.Service
	runs             *runsvc.Service
	files            *file.Service
	vault            *vault.Vault
	publisher        *events.Publisher
	logger           *slog.Logger
	publicURL        string
	now              func() time.Time
	httpClient       *http.Client
	feishuBaseURL    string
	feishuAccountURL string

	reconcileCh chan struct{}

	clientMu sync.Mutex
	clients  map[string]*cachedFeishuClient
}

type cachedFeishuClient struct {
	appID         string
	region        string
	secretVersion int
	client        *feishu.Client
}

// New constructs an integration Service.
func New(
	pool *pgxpool.Pool,
	agents *agent.Service,
	topics *topic.Service,
	runs *runsvc.Service,
	files *file.Service,
	publisher *events.Publisher,
	opts Options,
) *Service {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Service{
		pool:             pool,
		agents:           agents,
		topics:           topics,
		runs:             runs,
		files:            files,
		vault:            opts.Vault,
		publisher:        publisher,
		logger:           logger,
		publicURL:        strings.TrimRight(strings.TrimSpace(opts.PublicURL), "/"),
		now:              nowFn,
		httpClient:       opts.HTTPClient,
		feishuBaseURL:    strings.TrimRight(strings.TrimSpace(opts.FeishuBaseURL), "/"),
		feishuAccountURL: strings.TrimRight(strings.TrimSpace(opts.FeishuAccountURL), "/"),
		reconcileCh:      make(chan struct{}, 1),
		clients:          map[string]*cachedFeishuClient{},
	}
}

// Catalog returns the extensible list of integration providers.
func (s *Service) Catalog() []ProviderDescriptor {
	return DefaultCatalog()
}

// NotifyReconcile signals the background WebSocket manager to reconcile connections promptly.
func (s *Service) NotifyReconcile() {
	if s == nil || s.reconcileCh == nil {
		return
	}
	select {
	case s.reconcileCh <- struct{}{}:
	default:
	}
}

const integrationBaseColumns = `
	i.id::text, i.workspace_id::text, i.agent_id::text, coalesce(a.name, ''),
	i.provider, i.name, i.enabled, i.connection_mode, i.path_token, i.config,
	coalesce(i.secret_id::text, ''), i.secret_version, coalesce(i.delegated_by::text, ''),
	i.external_id, i.external_name, i.external_avatar, i.status, i.status_message,
	i.last_connected_at, i.last_event_at, i.last_error_at,
	i.inbound_count, i.outbound_count, coalesce(i.created_by::text, ''),
	i.version, i.created_at, i.updated_at`

const integrationColumns = integrationBaseColumns + `,
	(SELECT count(*) FROM agent_integration_threads th WHERE th.integration_id = i.id AND th.active = true)::int`

const integrationRuntimeColumns = integrationBaseColumns + `, 0::int`

type integrationRow struct {
	Integration
	PathToken string
	SecretID  string
}

type loadedIntegration struct {
	row     integrationRow
	secrets map[string]string
}

func scanIntegrationRow(row sqlkit.Scanner) (integrationRow, error) {
	var r integrationRow
	var cfgRaw []byte
	err := row.Scan(
		&r.ID, &r.WorkspaceID, &r.AgentID, &r.AgentName,
		&r.Provider, &r.Name, &r.Enabled, &r.ConnectionMode, &r.PathToken, &cfgRaw,
		&r.SecretID, &r.SecretVersion, &r.DelegatedBy,
		&r.ExternalID, &r.ExternalName, &r.ExternalAvatar, &r.Status, &r.StatusMessage,
		&r.LastConnectedAt, &r.LastEventAt, &r.LastErrorAt,
		&r.InboundCount, &r.OutboundCount, &r.CreatedBy,
		&r.Version, &r.CreatedAt, &r.UpdatedAt, &r.ThreadCount,
	)
	if err != nil {
		return integrationRow{}, err
	}
	r.Config = decodeAnyMap(cfgRaw)
	r.SecretConfigured = r.SecretID != "" && r.SecretVersion > 0
	r.LastConnectedAt = utcPtr(r.LastConnectedAt)
	r.LastEventAt = utcPtr(r.LastEventAt)
	r.LastErrorAt = utcPtr(r.LastErrorAt)
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return r, nil
}

func (s *Service) decorateIntegration(ctx context.Context, r integrationRow, includeCallback bool) Integration {
	var secrets map[string]string
	if r.SecretID != "" {
		if opened, err := s.openSecretMap(ctx, s.pool, r.WorkspaceID, r.SecretID, "agent_integration"); err == nil {
			secrets = opened
		}
	}
	return s.formatIntegration(r, secrets, includeCallback)
}

func (s *Service) decorateIntegrations(ctx context.Context, rows []integrationRow, includeCallback bool) []Integration {
	if len(rows) == 0 {
		return []Integration{}
	}
	secretIDs := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.SecretID != "" {
			secretIDs = append(secretIDs, r.SecretID)
		}
	}
	sealed := s.loadSealedSecretsByIDs(ctx, secretIDs, "agent_integration")
	out := make([]Integration, 0, len(rows))
	for _, r := range rows {
		secrets, _ := s.unsealRowSecret(r.WorkspaceID, r.SecretID, sealed)
		out = append(out, s.formatIntegration(r, secrets, includeCallback))
	}
	return out
}

func (s *Service) formatIntegration(r integrationRow, secrets map[string]string, includeCallback bool) Integration {
	out := r.Integration
	if len(secrets) > 0 {
		out.SecretFields = sortedKeys(secrets)
	}
	if includeCallback && r.PathToken != "" {
		out.CallbackPath = "/api/v1/integrations/" + r.Provider + "/events/" + r.PathToken
		if s.publicURL != "" {
			out.CallbackURL = s.publicURL + out.CallbackPath
		} else {
			out.CallbackURL = out.CallbackPath
		}
	}
	return out
}

// LoadAgentIntegrationSummaries batch-loads lightweight integration summaries for agent list/detail responses.
func (s *Service) LoadAgentIntegrationSummaries(ctx context.Context, workspaceID string, agents []agent.Agent) (map[string][]agent.IntegrationSummary, error) {
	if s == nil || s.pool == nil || len(agents) == 0 {
		return make(map[string][]agent.IntegrationSummary), nil
	}
	ids := make([]string, 0, len(agents))
	for _, item := range agents {
		ids = append(ids, item.ID)
	}
	return sqlkit.QueryGrouped(ctx, s.pool, `
		SELECT id::text, agent_id::text, provider, name, enabled, status, external_name
		FROM agent_integrations
		WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
		ORDER BY created_at ASC, id ASC`,
		func(sc sqlkit.Scanner) (string, agent.IntegrationSummary, error) {
			var agentID string
			var sum agent.IntegrationSummary
			err := sc.Scan(&sum.ID, &agentID, &sum.Provider, &sum.Name, &sum.Enabled, &sum.Status, &sum.ExternalName)
			return agentID, sum, err
		}, workspaceID, ids)
}

// ListForAgent lists all external integrations configured for an agent.
func (s *Service) ListForAgent(ctx context.Context, workspaceID, agentID string, actor Actor) ([]Integration, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor)
	if err != nil {
		return nil, err
	}
	rows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2
		ORDER BY i.created_at ASC, i.id ASC`, scanIntegrationRow, workspaceID, agentID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return s.decorateIntegrations(ctx, rows, s.isAgentManager(item, actor)), nil
}

// GetForAgent returns a single integration for an agent.
func (s *Service) GetForAgent(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor) (Integration, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor)
	if err != nil {
		return Integration{}, err
	}
	if _, err := uuid.Parse(integrationID); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	r, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.id = $3`,
		scanIntegrationRow, workspaceID, agentID, integrationID)
	if err != nil {
		return Integration{}, mapQueryError(err)
	}
	return s.decorateIntegration(ctx, r, s.isAgentManager(item, actor)), nil
}

// findByProviderAppID looks up an existing integration for the same agent, provider, and app_id.
func (s *Service) findByProviderAppID(ctx context.Context, workspaceID, agentID, provider, appID string, includeCallback bool) (Integration, bool, error) {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return Integration{}, false, nil
	}
	r, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.provider = $3 AND i.config->>'app_id' = $4
		ORDER BY i.created_at ASC, i.id ASC
		LIMIT 1`, scanIntegrationRow, workspaceID, agentID, provider, appID)
	if sqlkit.IsNotFound(err) {
		return Integration{}, false, nil
	}
	if err != nil {
		return Integration{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return s.decorateIntegration(ctx, r, includeCallback), true, nil
}

func (s *Service) loadAccessibleAgent(ctx context.Context, workspaceID, agentID string, actor Actor) (agent.Agent, error) {
	if s.agents == nil {
		return agent.Agent{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	viewerID := actor.UserID
	if viewerID == "" {
		viewerID = actor.ID
	}
	return s.agents.Get(ctx, workspaceID, agentID, viewerID, actor.ManagesAny)
}

func (s *Service) isAgentManager(item agent.Agent, actor Actor) bool {
	if actor.Kind == "agent" {
		return false
	}
	return actor.ManagesAny || (actor.UserID != "" && item.CreatedBy == actor.UserID)
}

func (s *Service) requireAgentManager(ctx context.Context, workspaceID, agentID string, actor Actor) (agent.Agent, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor)
	if err != nil {
		return agent.Agent{}, err
	}
	if !s.isAgentManager(item, actor) {
		return agent.Agent{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_manage_required"})
	}
	return item, nil
}

func (s *Service) requireWorkspaceMember(ctx context.Context, workspaceID, userID string) error {
	ok, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL)`,
		workspaceID, userID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if !ok {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "delegated_by", "reason": "member_not_found"})
	}
	return nil
}
