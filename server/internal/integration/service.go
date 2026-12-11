package integration

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"hash/fnv"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/file"
	runsvc "github.com/podgents/podgents/server/internal/run"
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

const integrationColumns = `
	i.id::text, i.workspace_id::text, i.agent_id::text, coalesce(a.name, ''),
	i.provider, i.name, i.enabled, i.connection_mode, i.path_token, i.config,
	coalesce(i.secret_id::text, ''), i.secret_version, coalesce(i.delegated_by::text, ''),
	i.external_id, i.external_name, i.external_avatar, i.status, i.status_message,
	i.last_connected_at, i.last_event_at, i.last_error_at,
	i.inbound_count, i.outbound_count, coalesce(i.created_by::text, ''),
	i.version, i.created_at, i.updated_at,
	(SELECT count(*) FROM agent_integration_threads th WHERE th.integration_id = i.id AND th.active = true)::int`

type integrationRow struct {
	Integration
	PathToken string
	SecretID  string
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanIntegrationRow(row rowScanner) (integrationRow, error) {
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
	out := r.Integration
	if r.SecretID != "" {
		if secrets, err := s.openSecretMap(ctx, s.pool, r.WorkspaceID, r.SecretID, "agent_integration"); err == nil {
			out.SecretFields = sortedKeys(secrets)
		}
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
	out := make(map[string][]agent.IntegrationSummary)
	if s == nil || s.pool == nil || len(agents) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(agents))
	for _, item := range agents {
		ids = append(ids, item.ID)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, agent_id::text, provider, name, enabled, status, external_name
		FROM agent_integrations
		WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
		ORDER BY created_at ASC, id ASC`, workspaceID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var agentID string
		var sum agent.IntegrationSummary
		if err := rows.Scan(&sum.ID, &agentID, &sum.Provider, &sum.Name, &sum.Enabled, &sum.Status, &sum.ExternalName); err != nil {
			return nil, err
		}
		out[agentID] = append(out[agentID], sum)
	}
	return out, rows.Err()
}

// ListForAgent lists all external integrations configured for an agent.
func (s *Service) ListForAgent(ctx context.Context, workspaceID, agentID string, actor Actor) ([]Integration, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor)
	if err != nil {
		return nil, err
	}
	isManager := s.isAgentManager(item, actor)
	rows, err := s.pool.Query(ctx, `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2
		ORDER BY i.created_at ASC, i.id ASC`, workspaceID, agentID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Integration, 0)
	for rows.Next() {
		r, err := scanIntegrationRow(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, s.decorateIntegration(ctx, r, isManager))
	}
	return out, rows.Err()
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
	r, err := scanIntegrationRow(s.pool.QueryRow(ctx, `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.id = $3`, workspaceID, agentID, integrationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Integration{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return s.decorateIntegration(ctx, r, s.isAgentManager(item, actor)), nil
}

// findByProviderAppID looks up an existing integration for the same agent, provider, and app_id.
func (s *Service) findByProviderAppID(ctx context.Context, workspaceID, agentID, provider, appID string, includeCallback bool) (Integration, bool, error) {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return Integration{}, false, nil
	}
	r, err := scanIntegrationRow(s.pool.QueryRow(ctx, `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.provider = $3 AND i.config->>'app_id' = $4
		ORDER BY i.created_at ASC, i.id ASC
		LIMIT 1`, workspaceID, agentID, provider, appID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Integration{}, false, nil
	}
	if err != nil {
		return Integration{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return s.decorateIntegration(ctx, r, includeCallback), true, nil
}

// integrationAppLockKey derives a deterministic PostgreSQL advisory lock key for one agent/provider/app tuple.
func integrationAppLockKey(workspaceID, agentID, provider, appID string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("agent_integration_app:"))
	_, _ = h.Write([]byte(workspaceID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(agentID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(provider))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(appID))
	return int64(h.Sum64())
}

// Create registers a new external integration for an agent, encrypts its secrets, and verifies connectivity.
func (s *Service) Create(ctx context.Context, workspaceID, agentID string, actor Actor, in CreateInput, meta RequestMeta) (Integration, error) {
	if s.vault == nil {
		return Integration{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	item, err := s.requireAgentManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return Integration{}, err
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider != ProviderFeishu {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "provider", "reason": "provider_unavailable"})
	}

	connMode := strings.ToLower(strings.TrimSpace(in.ConnectionMode))
	if connMode == "" {
		connMode = ConnModeWebSocket
	}
	if connMode != ConnModeWebSocket && connMode != ConnModeWebhook {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "connection_mode"})
	}

	cfg, err := normalizeFeishuConfig(in.Config)
	if err != nil {
		return Integration{}, err
	}
	secrets := cleanSecretMap(in.Secrets)
	if secrets["app_secret"] == "" {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "app_secret", "reason": "required"})
	}

	delegatedBy := strings.TrimSpace(in.DelegatedBy)
	if delegatedBy == "" {
		delegatedBy = actor.UserID
	}
	if delegatedBy == "" {
		delegatedBy = item.CreatedBy
	}
	if _, err := uuid.Parse(delegatedBy); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "delegated_by"})
	}
	if err := s.requireWorkspaceMember(ctx, workspaceID, delegatedBy); err != nil {
		return Integration{}, err
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	var botInfo feishu.BotInfo
	if !in.SkipVerify {
		client := s.newFeishuClient(stringVal(cfg, "app_id"), secrets["app_secret"], stringVal(cfg, "region"))
		info, verifyErr := client.GetBotInfo(ctx)
		if verifyErr != nil {
			return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field":  "app_secret",
				"reason": "feishu_credentials_invalid",
				"detail": verifyErr.Error(),
			})
		}
		botInfo = info
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		if botInfo.AppName != "" {
			name = botInfo.AppName
		} else {
			name = "飞书"
		}
	}
	if utf8.RuneCountInString(name) > MaxIntegrationNameRunes {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name", "reason": "too_long"})
	}

	pathToken, err := generatePathToken()
	if err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	initialStatus := StatusDisconnected
	if enabled {
		if connMode == ConnModeWebSocket {
			initialStatus = StatusConnecting
		} else {
			initialStatus = StatusConnected
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize concurrent creations for the same (workspace, agent, provider, app_id) and prevent duplicates.
	if appID := strings.TrimSpace(stringVal(cfg, "app_id")); appID != "" {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, integrationAppLockKey(workspaceID, agentID, provider, appID)); err != nil {
			return Integration{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		var existingID string
		err := tx.QueryRow(ctx, `
			SELECT id::text
			FROM agent_integrations
			WHERE workspace_id = $1 AND agent_id = $2 AND provider = $3 AND config->>'app_id' = $4
			ORDER BY created_at ASC, id ASC
			LIMIT 1`, workspaceID, agentID, provider, appID).Scan(&existingID)
		if err == nil {
			return Integration{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"field":          "app_id",
				"reason":         "integration_app_already_exists",
				"integration_id": existingID,
			})
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Integration{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
	}

	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM agent_integrations WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID).Scan(&count); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if count >= MaxIntegrationsPerAgent {
		return Integration{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "integration_limit_reached", "limit": MaxIntegrationsPerAgent})
	}

	secretID, err := s.storeSecretMapTx(ctx, tx, workspaceID, "agent_integration", provider+":"+name, secrets, 1)
	if err != nil {
		return Integration{}, err
	}
	cfgJSON, _ := json.Marshal(cfg)
	now := s.now().UTC()
	var createdBy any
	if _, parseErr := uuid.Parse(actor.UserID); parseErr == nil {
		createdBy = actor.UserID
	}

	var createdID string
	err = tx.QueryRow(ctx, `
		INSERT INTO agent_integrations (
			workspace_id, agent_id, provider, name, enabled, connection_mode, path_token,
			config, secret_id, secret_version, delegated_by,
			external_id, external_name, external_avatar, status, created_by, version, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::uuid,1,$10::uuid,$11,$12,$13,$14,$15,1,$16,$16)
		RETURNING id::text`,
		workspaceID, agentID, provider, name, enabled, connMode, pathToken,
		cfgJSON, secretID, delegatedBy,
		botInfo.OpenID, botInfo.AppName, botInfo.AvatarURL, initialStatus, createdBy, now).Scan(&createdID)
	if err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actor.Kind, ActorID: actor.ID,
		Action: "agent.integration.create", TargetKind: "agent", TargetID: agentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"integration_id": createdID, "provider": provider, "connection_mode": connMode, "enabled": enabled},
	}); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	created, err := s.GetForAgent(ctx, workspaceID, agentID, createdID, actor)
	if err != nil {
		return Integration{}, err
	}
	s.emitUpdated(ctx, workspaceID, actorEventSource(actor), created, "created", meta)
	s.NotifyReconcile()
	return created, nil
}

// Update partially updates an existing integration with optimistic concurrency checks.
func (s *Service) Update(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor, in UpdateInput, meta RequestMeta) (Integration, error) {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return Integration{}, err
	}
	if _, err := uuid.Parse(integrationID); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := scanIntegrationRow(tx.QueryRow(ctx, `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.id = $3
		FOR UPDATE OF i`, workspaceID, agentID, integrationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Integration{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if in.IfMatch != nil && *in.IfMatch != current.Version {
		return Integration{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": current.Version, "actual": *in.IfMatch,
		})
	}

	nextName := current.Name
	if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > MaxIntegrationNameRunes {
			return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
		}
		nextName = trimmed
	}
	nextEnabled := current.Enabled
	if in.Enabled != nil {
		nextEnabled = *in.Enabled
	}
	nextConnMode := current.ConnectionMode
	if in.ConnectionMode != nil {
		m := strings.ToLower(strings.TrimSpace(*in.ConnectionMode))
		if m != ConnModeWebSocket && m != ConnModeWebhook {
			return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "connection_mode"})
		}
		nextConnMode = m
	}
	nextDelegatedBy := current.DelegatedBy
	if in.DelegatedBy != nil && strings.TrimSpace(*in.DelegatedBy) != "" {
		d := strings.TrimSpace(*in.DelegatedBy)
		if _, err := uuid.Parse(d); err != nil {
			return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "delegated_by"})
		}
		if err := s.requireWorkspaceMember(ctx, workspaceID, d); err != nil {
			return Integration{}, err
		}
		nextDelegatedBy = d
	}

	mergedCfg := copyMap(current.Config)
	if in.Config != nil {
		for k, v := range in.Config {
			mergedCfg[k] = v
		}
	}
	nextCfg, err := normalizeFeishuConfig(mergedCfg)
	if err != nil {
		return Integration{}, err
	}

	// Prevent changing app_id to one already connected on another integration of the same agent.
	if nextAppID := strings.TrimSpace(stringVal(nextCfg, "app_id")); nextAppID != "" && nextAppID != strings.TrimSpace(stringVal(current.Config, "app_id")) {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, integrationAppLockKey(workspaceID, agentID, current.Provider, nextAppID)); err != nil {
			return Integration{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		var existingID string
		err := tx.QueryRow(ctx, `
			SELECT id::text
			FROM agent_integrations
			WHERE workspace_id = $1 AND agent_id = $2 AND provider = $3 AND config->>'app_id' = $4 AND id <> $5::uuid
			ORDER BY created_at ASC, id ASC
			LIMIT 1`, workspaceID, agentID, current.Provider, nextAppID, integrationID).Scan(&existingID)
		if err == nil {
			return Integration{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"field":          "app_id",
				"reason":         "integration_app_already_exists",
				"integration_id": existingID,
			})
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Integration{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
	}

	existingSecrets, err := s.openSecretMap(ctx, tx, workspaceID, current.SecretID, "agent_integration")
	if err != nil {
		existingSecrets = map[string]string{}
	}
	secretsChanged := false
	switch strings.ToLower(strings.TrimSpace(in.SecretOperation)) {
	case "clear":
		existingSecrets = map[string]string{}
		secretsChanged = true
	default:
		for _, k := range in.ClearSecrets {
			tk := strings.TrimSpace(k)
			if _, ok := existingSecrets[tk]; ok {
				delete(existingSecrets, tk)
				secretsChanged = true
			}
		}
		for k, v := range cleanSecretMap(in.Secrets) {
			if existingSecrets[k] != v {
				existingSecrets[k] = v
				secretsChanged = true
			}
		}
	}
	if existingSecrets["app_secret"] == "" {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "app_secret", "reason": "required"})
	}

	extID, extName, extAvatar := current.ExternalID, current.ExternalName, current.ExternalAvatar
	credsChanged := secretsChanged || stringVal(nextCfg, "app_id") != stringVal(current.Config, "app_id") || stringVal(nextCfg, "region") != stringVal(current.Config, "region")
	if credsChanged && !in.SkipVerify {
		client := s.newFeishuClient(stringVal(nextCfg, "app_id"), existingSecrets["app_secret"], stringVal(nextCfg, "region"))
		info, verifyErr := client.GetBotInfo(ctx)
		if verifyErr != nil {
			return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field":  "app_secret",
				"reason": "feishu_credentials_invalid",
				"detail": verifyErr.Error(),
			})
		}
		extID, extName, extAvatar = info.OpenID, info.AppName, info.AvatarURL
	}

	nextSecretID := current.SecretID
	nextSecretVersion := current.SecretVersion
	now := s.now().UTC()
	if secretsChanged {
		nextSecretVersion = current.SecretVersion + 1
		newID, err := s.storeSecretMapTx(ctx, tx, workspaceID, "agent_integration", current.Provider+":"+nextName, existingSecrets, nextSecretVersion)
		if err != nil {
			return Integration{}, err
		}
		if current.SecretID != "" {
			_, _ = tx.Exec(ctx, `UPDATE secrets SET cleared_at = $3, updated_at = $3 WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`,
				workspaceID, current.SecretID, now)
		}
		nextSecretID = newID
	}

	nextStatus := current.Status
	nextStatusMsg := current.StatusMessage
	if !nextEnabled {
		nextStatus = StatusDisconnected
		nextStatusMsg = ""
	} else if nextConnMode == ConnModeWebhook {
		nextStatus = StatusConnected
		nextStatusMsg = ""
	} else if !current.Enabled || current.ConnectionMode != ConnModeWebSocket || credsChanged {
		nextStatus = StatusConnecting
		nextStatusMsg = ""
	}

	cfgJSON, _ := json.Marshal(nextCfg)
	if _, err := tx.Exec(ctx, `
		UPDATE agent_integrations
		SET name = $4, enabled = $5, connection_mode = $6, config = $7,
		    secret_id = NULLIF($8,'')::uuid, secret_version = $9,
		    delegated_by = NULLIF($10,'')::uuid,
		    external_id = $11, external_name = $12, external_avatar = $13,
		    status = $14, status_message = $15,
		    version = version + 1, updated_at = $16
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		workspaceID, agentID, integrationID,
		nextName, nextEnabled, nextConnMode, cfgJSON,
		nextSecretID, nextSecretVersion, nextDelegatedBy,
		extID, extName, extAvatar, nextStatus, nextStatusMsg, now); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actor.Kind, ActorID: actor.ID,
		Action: "agent.integration.update", TargetKind: "agent", TargetID: agentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"integration_id": integrationID, "enabled": nextEnabled, "connection_mode": nextConnMode},
	}); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.dropCachedClient(integrationID)
	updated, err := s.GetForAgent(ctx, workspaceID, agentID, integrationID, actor)
	if err != nil {
		return Integration{}, err
	}
	s.emitUpdated(ctx, workspaceID, actorEventSource(actor), updated, "updated", meta)
	s.NotifyReconcile()
	return updated, nil
}

// Delete removes an integration, clears its encrypted secret, and stops any live transport.
func (s *Service) Delete(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor, meta RequestMeta) error {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return err
	}
	if _, err := uuid.Parse(integrationID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var provider, secretID string
	err = tx.QueryRow(ctx, `
		DELETE FROM agent_integrations
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING provider, coalesce(secret_id::text, '')`,
		workspaceID, agentID, integrationID).Scan(&provider, &secretID)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	now := s.now().UTC()
	if secretID != "" {
		_, _ = tx.Exec(ctx, `UPDATE secrets SET cleared_at = $3, updated_at = $3 WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`,
			workspaceID, secretID, now)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actor.Kind, ActorID: actor.ID,
		Action: "agent.integration.delete", TargetKind: "agent", TargetID: agentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"integration_id": integrationID, "provider": provider},
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.dropCachedClient(integrationID)
	s.emitUpdated(ctx, workspaceID, actorEventSource(actor), Integration{
		ID: integrationID, WorkspaceID: workspaceID, AgentID: agentID, Provider: provider,
	}, "deleted", meta)
	s.NotifyReconcile()
	return nil
}

// TestConnection verifies credentials against Feishu and optionally delivers a test card.
func (s *Service) TestConnection(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor, in TestInput) (TestResult, error) {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return TestResult{}, err
	}
	row, secrets, err := s.loadIntegrationWithSecrets(ctx, workspaceID, agentID, integrationID)
	if err != nil {
		return TestResult{}, err
	}
	if row.Provider != ProviderFeishu {
		return TestResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "provider_unavailable"})
	}
	client := s.newFeishuClient(stringVal(row.Config, "app_id"), secrets["app_secret"], stringVal(row.Config, "region"))
	info, err := client.GetBotInfo(ctx)
	if err != nil {
		return TestResult{OK: false, Detail: err.Error()}, nil
	}
	// Refresh bot identity metadata on successful test.
	_, _ = s.pool.Exec(ctx, `
		UPDATE agent_integrations
		SET external_id = $3, external_name = $4, external_avatar = $5, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, integrationID, info.OpenID, info.AppName, info.AvatarURL)

	res := TestResult{
		OK:             true,
		ExternalID:     info.OpenID,
		ExternalName:   info.AppName,
		ExternalAvatar: info.AvatarURL,
	}

	receiveID := strings.TrimSpace(in.ReceiveID)
	receiveType := strings.TrimSpace(in.ReceiveIDType)
	if receiveID == "" && actor.UserID != "" {
		// If the caller bound their own Feishu account, send a quick verification DM to them when requested with text.
		if strings.TrimSpace(in.Text) != "" {
			if bound, ok := s.findExternalIdentityByUser(ctx, workspaceID, actor.UserID, ProviderFeishu); ok {
				receiveID = bound.ExternalUserID
				receiveType = "open_id"
			}
		}
	}
	if receiveID != "" {
		if receiveType == "" {
			receiveType = "chat_id"
		}
		text := strings.TrimSpace(in.Text)
		if text == "" {
			text = "PodGents 连接测试成功，智能体 **" + row.AgentName + "** 已就绪。"
		}
		card := feishu.BuildAgentReplyCard(row.AgentName, text, "")
		msgID, sendErr := client.SendMessage(ctx, receiveType, receiveID, "interactive", feishu.CardJSON(card))
		if sendErr != nil {
			res.OK = false
			res.Detail = sendErr.Error()
			return res, nil
		}
		res.MessageID = msgID
	}
	return res, nil
}

// Reconnect forces the WebSocket manager to re-establish the integration's long connection.
func (s *Service) Reconnect(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor) error {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return err
	}
	if _, err := uuid.Parse(integrationID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE agent_integrations
		SET version = version + 1, status = CASE WHEN enabled AND connection_mode = 'websocket' THEN 'connecting' ELSE status END, status_message = '', updated_at = now()
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`, workspaceID, agentID, integrationID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	s.dropCachedClient(integrationID)
	s.NotifyReconcile()
	return nil
}

// SendMessage proactively pushes a message or interactive card through an agent's Feishu integration.
// Usable by managers or by the agent itself during an active run.
func (s *Service) SendMessage(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor, in SendInput) (SendResult, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor); err != nil {
		return SendResult{}, err
	}
	if actor.Kind == "agent" && actor.ID != agentID {
		return SendResult{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "integration_agent_mismatch"})
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return SendResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "text", "reason": "required"})
	}
	row, secrets, err := s.loadIntegrationWithSecrets(ctx, workspaceID, agentID, integrationID)
	if err != nil {
		return SendResult{}, err
	}
	if !row.Enabled {
		return SendResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "integration_disabled"})
	}
	if row.Provider != ProviderFeishu {
		return SendResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "provider_unavailable"})
	}

	receiveType := strings.TrimSpace(in.ReceiveIDType)
	receiveID := strings.TrimSpace(in.ReceiveID)
	if receiveID == "" {
		// Fall back to the most recently active chat bound to this integration.
		var latestChatID string
		_ = s.pool.QueryRow(ctx, `
			SELECT external_chat_id FROM agent_integration_threads
			WHERE integration_id = $1 AND active = true
			ORDER BY last_activity_at DESC LIMIT 1`, integrationID).Scan(&latestChatID)
		if latestChatID != "" {
			receiveType = "chat_id"
			receiveID = latestChatID
		} else if actor.UserID != "" {
			if bound, ok := s.findExternalIdentityByUser(ctx, workspaceID, actor.UserID, ProviderFeishu); ok {
				receiveType = "open_id"
				receiveID = bound.ExternalUserID
			}
		}
	}
	if receiveID == "" {
		return SendResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "receive_id", "reason": "required"})
	}
	if receiveType == "" {
		receiveType = "chat_id"
	}

	client := s.clientForRow(row, secrets)
	format := strings.ToLower(strings.TrimSpace(in.Format))
	if format == "" {
		format = ReplyFormatCard
	}
	var msgID string
	if format == ReplyFormatText {
		msgID, err = client.SendMessage(ctx, receiveType, receiveID, "text", feishu.TextContentJSON(text))
	} else {
		title := strings.TrimSpace(in.Title)
		if title == "" {
			title = row.AgentName
		}
		linkURL := s.resolveDeepLink(in.Link)
		var card map[string]any
		if linkURL != "" {
			card = feishu.BuildNotificationCard("info", title, text, linkURL, "")
		} else {
			card = feishu.BuildAgentReplyCard(title, text, "")
		}
		msgID, err = client.SendMessage(ctx, receiveType, receiveID, "interactive", feishu.CardJSON(card))
	}
	if err != nil {
		return SendResult{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "feishu_delivery_failed", "detail": err.Error()})
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE agent_integrations SET outbound_count = outbound_count + 1, updated_at = now()
		WHERE id = $1`, integrationID)
	return SendResult{MessageID: msgID, ReceiveIDType: receiveType, ReceiveID: receiveID}, nil
}

// ListThreads returns active external chat/thread to PodGents topic mappings for an integration.
func (s *Service) ListThreads(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor) ([]ThreadBinding, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(integrationID); err != nil {
		return nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT th.id::text, th.integration_id::text, th.agent_id::text,
		       th.external_chat_id, th.external_thread_key, th.chat_type, th.chat_name,
		       th.topic_id::text, coalesce(t.title, ''), th.last_external_message_id,
		       th.last_activity_at, th.active, th.created_at
		FROM agent_integration_threads th
		LEFT JOIN topics t ON t.id = th.topic_id AND t.workspace_id = th.workspace_id
		WHERE th.workspace_id = $1 AND th.agent_id = $2 AND th.integration_id = $3 AND th.active = true
		ORDER BY th.last_activity_at DESC
		LIMIT 50`, workspaceID, agentID, integrationID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]ThreadBinding, 0)
	for rows.Next() {
		var item ThreadBinding
		if err := rows.Scan(
			&item.ID, &item.IntegrationID, &item.AgentID,
			&item.ExternalChatID, &item.ExternalThreadKey, &item.ChatType, &item.ChatName,
			&item.TopicID, &item.TopicTitle, &item.LastExternalMessageID,
			&item.LastActivityAt, &item.Active, &item.CreatedAt,
		); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.LastActivityAt = item.LastActivityAt.UTC()
		item.CreatedAt = item.CreatedAt.UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// UnbindThread deactivates one chat-to-topic thread mapping so the next message opens a fresh topic.
func (s *Service) UnbindThread(ctx context.Context, workspaceID, agentID, integrationID, threadID string, actor Actor) error {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return err
	}
	if _, err := uuid.Parse(threadID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE agent_integration_threads
		SET active = false, updated_at = now()
		WHERE workspace_id = $1 AND agent_id = $2 AND integration_id = $3 AND id = $4 AND active = true`,
		workspaceID, agentID, integrationID, threadID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if row, secrets, loadErr := s.loadIntegrationByID(ctx, integrationID); loadErr == nil && row.Provider == ProviderFeishu {
		s.clearThreadPendingReactions(ctx, threadID, s.clientForRow(row, secrets))
	}
	return nil
}

// --- Helpers ---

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
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL)`,
		workspaceID, userID).Scan(&ok)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if !ok {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "delegated_by", "reason": "member_not_found"})
	}
	return nil
}

func (s *Service) loadIntegrationWithSecrets(ctx context.Context, workspaceID, agentID, integrationID string) (integrationRow, map[string]string, error) {
	if _, err := uuid.Parse(integrationID); err != nil {
		return integrationRow{}, nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	row, err := scanIntegrationRow(s.pool.QueryRow(ctx, `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.id = $3`, workspaceID, agentID, integrationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return integrationRow{}, nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return integrationRow{}, nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	secrets, err := s.openSecretMap(ctx, s.pool, workspaceID, row.SecretID, "agent_integration")
	if err != nil {
		return integrationRow{}, nil, err
	}
	return row, secrets, nil
}

func (s *Service) loadIntegrationByPathToken(ctx context.Context, provider, pathToken string) (integrationRow, map[string]string, error) {
	row, err := scanIntegrationRow(s.pool.QueryRow(ctx, `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
		WHERE i.provider = $1 AND i.path_token = $2`, provider, strings.TrimSpace(pathToken)))
	if errors.Is(err, pgx.ErrNoRows) {
		return integrationRow{}, nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return integrationRow{}, nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	secrets, err := s.openSecretMap(ctx, s.pool, row.WorkspaceID, row.SecretID, "agent_integration")
	if err != nil {
		return integrationRow{}, nil, err
	}
	return row, secrets, nil
}

func (s *Service) loadIntegrationByID(ctx context.Context, integrationID string) (integrationRow, map[string]string, error) {
	row, err := scanIntegrationRow(s.pool.QueryRow(ctx, `
		SELECT `+integrationColumns+`
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
		WHERE i.id = $1`, integrationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return integrationRow{}, nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return integrationRow{}, nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	secrets, err := s.openSecretMap(ctx, s.pool, row.WorkspaceID, row.SecretID, "agent_integration")
	if err != nil {
		return integrationRow{}, nil, err
	}
	return row, secrets, nil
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

func (s *Service) storeSecretMapTx(ctx context.Context, tx pgx.Tx, workspaceID, purpose, hint string, secrets map[string]string, secretVersion int) (string, error) {
	if s.vault == nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	raw, err := json.Marshal(secrets)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	sealed, err := s.vault.Seal(raw)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	var secretID string
	err = tx.QueryRow(ctx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id::text`,
		workspaceID, purpose, truncateRunes(hint, 96), sealed, s.vault.Version(), secretVersion).Scan(&secretID)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	return secretID, nil
}

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Service) openSecretMap(ctx context.Context, q queryRower, workspaceID, secretID, purpose string) (map[string]string, error) {
	if secretID == "" || s.vault == nil {
		return map[string]string{}, nil
	}
	var ciphertext []byte
	err := q.QueryRow(ctx, `
		SELECT ciphertext FROM secrets
		WHERE workspace_id = $1 AND id = $2 AND purpose = $3 AND cleared_at IS NULL`,
		workspaceID, secretID, purpose).Scan(&ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	plain, err := s.vault.Open(ciphertext)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	var out map[string]string
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}

func (s *Service) emitUpdated(ctx context.Context, workspaceID string, source v1.EventSource, item Integration, action string, meta RequestMeta) {
	if s.publisher == nil {
		return
	}
	payload, err := json.Marshal(v1.AgentIntegrationUpdatedPayload{
		IntegrationID: item.ID,
		Provider:      item.Provider,
		Action:        action,
		Status:        item.Status,
		Enabled:       item.Enabled,
		Version:       item.Version,
	})
	if err != nil {
		return
	}
	traceID := strings.TrimSpace(meta.TraceID)
	if traceID == "" {
		traceID = strings.TrimSpace(meta.RequestID)
	}
	if traceID == "" {
		traceID = uuid.NewString()
	}
	_, _ = s.publisher.Append(ctx, v1.EventEnvelope{
		EventID:       uuid.NewString(),
		Type:          v1.EventAgentIntegrationUpdated,
		SchemaVersion: v1.SchemaVersion,
		WorkspaceID:   workspaceID,
		OccurredAt:    s.now().UTC(),
		Source:        source,
		Subject:       v1.Subject{AgentID: item.AgentID},
		Causality:     v1.Causality{TraceID: traceID},
		Payload:       payload,
	})
}

func (s *Service) topicURL(topicID string) string {
	if s.publicURL == "" || strings.TrimSpace(topicID) == "" {
		return ""
	}
	return s.publicURL + "/#/topics/" + strings.TrimSpace(topicID)
}

func (s *Service) resolveDeepLink(link string) string {
	trimmed := strings.TrimSpace(link)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://") {
		return trimmed
	}
	if s.publicURL == "" {
		return ""
	}
	rel := strings.TrimLeft(trimmed, "/")
	rel = strings.TrimPrefix(rel, "#/")
	rel = strings.TrimPrefix(rel, "#")
	rel = strings.TrimLeft(rel, "/")
	if rel == "" {
		return s.publicURL
	}
	return s.publicURL + "/#/" + rel
}

func normalizeFeishuConfig(raw map[string]any) (map[string]any, error) {
	appID := strings.TrimSpace(stringVal(raw, "app_id"))
	if appID == "" || len(appID) > 128 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "app_id", "reason": "required"})
	}
	region := feishu.NormalizeRegion(stringVal(raw, "region"))

	sessionMode := strings.ToLower(strings.TrimSpace(stringVal(raw, "session_mode")))
	if sessionMode == "" {
		sessionMode = SessionModePerChat
	}
	if sessionMode != SessionModePerChat && sessionMode != SessionModeBotHome {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "session_mode"})
	}

	groupPolicy := strings.ToLower(strings.TrimSpace(stringVal(raw, "group_policy")))
	if groupPolicy == "" {
		groupPolicy = GroupPolicyMentionOnly
	}
	if groupPolicy != GroupPolicyMentionOnly && groupPolicy != GroupPolicyAll {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "group_policy"})
	}

	replyFormat := strings.ToLower(strings.TrimSpace(stringVal(raw, "reply_format")))
	if replyFormat == "" {
		replyFormat = ReplyFormatCard
	}
	if replyFormat != ReplyFormatCard && replyFormat != ReplyFormatText {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "reply_format"})
	}

	identityMode := strings.ToLower(strings.TrimSpace(stringVal(raw, "identity_mode")))
	if identityMode == "" {
		identityMode = IdentityModeDelegatedFallback
	}
	if identityMode != IdentityModeDelegatedFallback && identityMode != IdentityModeBoundOnly {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "identity_mode"})
	}

	replyInThread := boolVal(raw, "reply_in_thread", true)
	interactiveApprovals := boolVal(raw, "interactive_approvals", true)
	reactionAck := boolVal(raw, "reaction_ack", true)
	allowedChatIDs := stringSliceVal(raw, "allowed_chat_ids")

	return map[string]any{
		"region":                region,
		"app_id":                appID,
		"session_mode":          sessionMode,
		"group_policy":          groupPolicy,
		"reply_format":          replyFormat,
		"reply_in_thread":       replyInThread,
		"identity_mode":         identityMode,
		"interactive_approvals": interactiveApprovals,
		"reaction_ack":          reactionAck,
		"allowed_chat_ids":      allowedChatIDs,
	}, nil
}

func generatePathToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return PathTokenPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

func actorEventSource(a Actor) v1.EventSource {
	switch a.Kind {
	case "user":
		return v1.EventSource{Kind: v1.SourceKindUser, ID: a.ID}
	case "agent":
		return v1.EventSource{Kind: v1.SourceKindAgent, ID: a.ID}
	default:
		return v1.EventSource{Kind: v1.SourceKindSystem, ID: "integration"}
	}
}

func cleanSecretMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		tk := strings.TrimSpace(k)
		tv := strings.TrimSpace(v)
		if tk != "" && tv != "" {
			out[tk] = tv
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		if strings.TrimSpace(v) != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func decodeAnyMap(raw []byte) map[string]any {
	out := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out
}

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func stringVal(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func boolVal(m map[string]any, key string, fallback bool) bool {
	if m == nil {
		return fallback
	}
	if b, ok := m[key].(bool); ok {
		return b
	}
	return fallback
}

func stringSliceVal(m map[string]any, key string) []string {
	if m == nil {
		return []string{}
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return []string{}
	}
	out := []string{}
	seen := map[string]bool{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	switch list := raw.(type) {
	case []string:
		for _, item := range list {
			add(item)
		}
	case []any:
		for _, item := range list {
			if s, ok := item.(string); ok {
				add(s)
			}
		}
	}
	return out
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}
